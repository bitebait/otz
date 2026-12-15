// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bitebait/otz/internal/tools"
)

func TestXMLLoaderCachesEachPathPerReload(t *testing.T) {
	doc := &tools.XMLDoc{Root: &tools.XMLNode{Name: "monster"}}
	readErr := errors.New("missing monster")
	reads := map[string]int{}
	read := func(path string) (*tools.XMLDoc, error) {
		reads[path]++
		if path == "missing.xml" {
			return nil, readErr
		}
		return doc, nil
	}
	cached := CacheXMLLoader(read)
	cases := []struct {
		name    string
		path    string
		wantDoc *tools.XMLDoc
		wantErr error
	}{
		{name: "document", path: "monster.xml", wantDoc: doc},
		{name: "error", path: "missing.xml", wantErr: readErr},
	}

	t.Run("concurrent reads", func(t *testing.T) {
		for range 4 {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					got, err := cached.Read(tc.path)
					if got != tc.wantDoc {
						t.Errorf("document for %q = %v, want %v", tc.path, got, tc.wantDoc)
					}
					if err != tc.wantErr {
						t.Errorf("error for %q = %v, want %v", tc.path, err, tc.wantErr)
					}
				})
			}
		}
	})
	if reads["monster.xml"] != 1 || reads["missing.xml"] != 1 {
		t.Fatalf("backing reads = %v, want one per path", reads)
	}

	next := CacheXMLLoader(read)
	if got, err := next.Read("monster.xml"); got != doc || err != nil || reads["monster.xml"] != 2 {
		t.Errorf("new reload: document = %v, error = %v, reads = %v", got, err, reads)
	}
}

func TestPrepareMonsterReloadXMLReplaysReads(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "monsters.xml")
	shared := filepath.Join(dir, "shared.xml")
	missing := filepath.Join(dir, "missing.xml")
	broken := filepath.Join(dir, "broken.xml")
	sources := map[string]string{
		index: `<monsters>
			<!-- Entries without both attributes are ignored. -->
			<other name="Other" file="ignored.xml"/>
			<monster name="NoFile"/>
			<monster file="ignored.xml"/>
			<monster name="A" file="shared.xml"/>
			<monster name="Missing A" file="missing.xml"/>
			<monster name="Broken" file="broken.xml"/>
			<monster name="Missing B" file="missing.xml"/>
			<monster name="B" file="shared.xml"/>
		</monsters>`,
		shared: `<monster name="Shared"><health now="5" max="6"/></monster>`,
		broken: `<monster`,
	}
	read := func(path string) (*tools.XMLDoc, error) {
		source, ok := sources[path]
		if !ok {
			return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
		}
		return tools.ParseXML(path, []byte(source))
	}

	base, wantWarnings, err := LoadMonstersWith(index, nil, MonsterOptions{ReadXML: read})
	if err != nil || base.Len() != 2 || len(wantWarnings) != 7 {
		t.Fatalf("direct load: catalog = %v, warnings = %v, error = %v", base, wantWarnings, err)
	}

	var calls []string
	countReads := func(path string) (*tools.XMLDoc, error) {
		calls = append(calls, path)
		return read(path)
	}
	ctx := t.Context()
	prepared, err := PrepareMonsterReloadXML(ctx, index, countReads)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{index, shared, missing, broken}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("preparation reads = %v, want %v", calls, wantCalls)
	}

	sources[shared] = `<monster name="Edited"><health now="9" max="9"/></monster>`
	sources[missing] = sources[shared]
	loaded, warnings, err := LoadMonstersWith(index, nil, MonsterOptions{ReadXML: prepared})
	if err != nil || loaded.Len() != 2 || !slices.Equal(warnings, wantWarnings) {
		t.Fatalf("prepared load: catalog = %v, warnings = %v, error = %v", loaded, warnings, err)
	}
	for _, name := range []string{"A", "B"} {
		got, want := loaded.Get(name), base.Get(name)
		if got == nil || got.ID != want.ID || got.Name != want.Name || got.Health != want.Health || got.HealthMax != want.HealthMax {
			t.Errorf("prepared %s = %+v, want %+v", name, got, want)
		}
	}
	if doc, err := prepared.Read(filepath.Join(dir, "ignored.xml")); doc != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("unprepared path: document = %v, error = %v", doc, err)
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("backing reads after reuse = %v, want %v", calls, wantCalls)
	}

	next, err := PrepareMonsterReloadXML(ctx, index, read)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, warnings, err := loaded.Reload(index, nil, MonsterOptions{ReadXML: next})
	if err != nil || reloaded.Len() != 4 || len(warnings) != 3 {
		t.Fatalf("next reload: catalog = %v, warnings = %v, error = %v", reloaded, warnings, err)
	}
	if got := reloaded.Get("A"); got == nil || got.ID != loaded.Get("A").ID || got.Name != "Edited" || got.Health != 9 {
		t.Errorf("reloaded monster = %+v", got)
	}
}

func TestPrepareMonsterReloadXMLReappliesSpells(t *testing.T) {
	reads := 0
	read := func(path string) (*tools.XMLDoc, error) {
		reads++
		body := `<monster name="A"><health now="5" max="6"/><attacks><attack name="custom"/></attacks></monster>`
		if path == "monsters.xml" {
			body = `<monsters><monster name="A" file="a.xml"/></monsters>`
		}
		return tools.ParseXML(path, []byte(body))
	}

	prepared, err := PrepareMonsterReloadXML(t.Context(), "monsters.xml", read)
	if err != nil {
		t.Fatal(err)
	}
	opts := MonsterOptions{ReadXML: prepared}
	first, warnings, err := LoadMonstersWith("monsters.xml", nil, opts)
	if err != nil || len(warnings) != 2 {
		t.Fatalf("first load: warnings = %v, error = %v", warnings, err)
	}
	if a := first.Get("A"); a == nil || len(a.Attacks) != 0 {
		t.Fatalf("first load: monster = %+v", a)
	}

	opts.SpellExists = func(name string) bool { return name == "custom" }
	second, warnings, err := first.Reload("monsters.xml", nil, opts)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("second load: warnings = %v, error = %v", warnings, err)
	}
	if a := second.Get("A"); a == nil || len(a.Attacks) != 1 || a.Attacks[0].Kind != MonsterSpellRegistered {
		t.Errorf("second load: monster = %+v", a)
	}
	if reads != 2 || len(first.Get("A").Attacks) != 0 {
		t.Errorf("XML reads = %d, original attacks = %v", reads, first.Get("A").Attacks)
	}
}

func TestPrepareMonsterReloadXMLIndexFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		readErr    error
	}{
		{name: "missing", readErr: fs.ErrNotExist},
		{name: "parse error", body: `<monsters><monster`},
		{name: "wrong root", body: `<other><monster name="A" file="a.xml"/></other>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(path string) (*tools.XMLDoc, error) {
				if path != "monsters.xml" {
					t.Fatalf("read definition %q with an invalid index", path)
				}
				if tc.readErr != nil {
					return nil, tc.readErr
				}
				return tools.ParseXML(path, []byte(tc.body))
			}
			prepared, err := PrepareMonsterReloadXML(t.Context(), "monsters.xml", read)
			if prepared != nil || err == nil {
				t.Fatalf("invalid index: has loader = %t, error = %v", prepared != nil, err)
			}
			if tc.readErr != nil && !errors.Is(err, tc.readErr) {
				t.Errorf("error = %v, want %v", err, tc.readErr)
			}
		})
	}
}

func TestPrepareMonsterReloadXMLCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, cancelOn string
		wantCalls      []string
	}{
		{name: "before reading"},
		{name: "during index", cancelOn: "monsters.xml", wantCalls: []string{"monsters.xml"}},
		{name: "during definition", cancelOn: "a.xml", wantCalls: []string{"monsters.xml", "a.xml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelOn == "" {
				cancel()
			}
			var calls []string
			read := func(path string) (*tools.XMLDoc, error) {
				calls = append(calls, path)
				if path == tc.cancelOn {
					cancel()
				}
				if path == "monsters.xml" {
					return tools.ParseXML(path, []byte(`<monsters><monster name="A" file="a.xml"/><monster name="B" file="b.xml"/></monsters>`))
				}
				return tools.ParseXML(path, []byte(`<monster name="A"><health now="5" max="6"/></monster>`))
			}
			prepared, err := PrepareMonsterReloadXML(ctx, "monsters.xml", read)
			if prepared != nil || !errors.Is(err, context.Canceled) || !slices.Equal(calls, tc.wantCalls) {
				t.Errorf("canceled: has loader = %t, error = %v, calls = %v", prepared != nil, err, calls)
			}
		})
	}
}

func TestXMLLoaderCleansCacheKeysAndPreservesRawPath(t *testing.T) {
	dir := t.TempDir()
	cleanDoc := filepath.Join(dir, "monster.xml")
	cleanErr := filepath.Join(dir, "missing.xml")
	cleanOther := filepath.Join(dir, "other", "monster.xml")

	rawDocFirst := dir + string(filepath.Separator) + "sub/../monster.xml"
	rawErrFirst := dir + "/./missing.xml"
	rawOther := dir + "/other/./monster.xml"

	docMain := &tools.XMLDoc{Root: &tools.XMLNode{Name: "monster"}}
	docOther := &tools.XMLDoc{Root: &tools.XMLNode{Name: "other"}}
	readErr := errors.New("missing monster")

	var rawCalls []string
	read := func(path string) (*tools.XMLDoc, error) {
		rawCalls = append(rawCalls, path)
		switch filepath.Clean(path) {
		case cleanDoc:
			return docMain, nil
		case cleanOther:
			return docOther, nil
		default:
			return nil, readErr
		}
	}
	cached := CacheXMLLoader(read)

	cases := []struct {
		name      string
		path      string
		wantDoc   *tools.XMLDoc
		wantErr   error
		wantCalls []string
	}{
		{
			name:      "seed raw document path",
			path:      rawDocFirst,
			wantDoc:   docMain,
			wantCalls: []string{rawDocFirst},
		},
		{
			name:      "clean document path hits cache",
			path:      cleanDoc,
			wantDoc:   docMain,
			wantCalls: []string{rawDocFirst},
		},
		{
			name:      "duplicate slash document path hits cache",
			path:      dir + "//monster.xml",
			wantDoc:   docMain,
			wantCalls: []string{rawDocFirst},
		},
		{
			name:      "seed raw error path",
			path:      rawErrFirst,
			wantErr:   readErr,
			wantCalls: []string{rawDocFirst, rawErrFirst},
		},
		{
			name:      "clean error path hits cache",
			path:      cleanErr,
			wantErr:   readErr,
			wantCalls: []string{rawDocFirst, rawErrFirst},
		},
		{
			name:      "distinct cleaned path misses cache",
			path:      rawOther,
			wantDoc:   docOther,
			wantCalls: []string{rawDocFirst, rawErrFirst, rawOther},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cached.Read(tc.path)
			if got != tc.wantDoc {
				t.Errorf("document for %q = %v, want %v", tc.path, got, tc.wantDoc)
			}
			if err != tc.wantErr {
				t.Errorf("error for %q = %v, want %v", tc.path, err, tc.wantErr)
			}
			if !slices.Equal(rawCalls, tc.wantCalls) {
				t.Errorf("backing reads = %v, want %v", rawCalls, tc.wantCalls)
			}
		})
	}
}

func TestPrepareMonsterReloadXMLCleansCacheKeys(t *testing.T) {
	dir := t.TempDir()
	cleanIndex := filepath.Join(dir, "monster", "monsters.xml")
	cleanDef := filepath.Join(dir, "monster", "nested", "a.xml")
	prepareIndex := dir + string(filepath.Separator) + "monster/./monsters.xml"
	splitDir, _ := filepath.Split(prepareIndex)
	wantRawDef := splitDir + "nested/./a.xml"

	sources := map[string]string{
		cleanIndex: `<monsters>
			<monster name="A" file="nested/./a.xml"/>
			<monster name="B" file="nested/sub/../a.xml"/>
		</monsters>`,
		cleanDef: `<monster name="Shared"><health now="5" max="6"/></monster>`,
	}

	var rawCalls []string
	read := func(path string) (*tools.XMLDoc, error) {
		rawCalls = append(rawCalls, path)
		body, ok := sources[filepath.Clean(path)]
		if !ok {
			return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrNotExist}
		}
		return tools.ParseXML(path, []byte(body))
	}

	prepared, err := PrepareMonsterReloadXML(t.Context(), prepareIndex, read)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{prepareIndex, wantRawDef}
	if !slices.Equal(rawCalls, wantCalls) {
		t.Fatalf("preparation reads = %v, want %v", rawCalls, wantCalls)
	}

	loaded, warnings, err := LoadMonstersWith(cleanIndex, nil, MonsterOptions{ReadXML: prepared})
	if err != nil || len(warnings) != 0 || loaded.Len() != 2 {
		t.Fatalf("prepared load: len = %d, warnings = %v, error = %v", loaded.Len(), warnings, err)
	}

	missCases := []struct {
		name string
		path string
	}{
		{name: "uncleaned sibling path", path: dir + string(filepath.Separator) + "monster/./other.xml"},
		{name: "parent directory basename collision", path: dir + "/monster/nested/../a.xml"},
		{name: "separate directory same filename", path: filepath.Join(dir, "other", "a.xml")},
	}
	for _, tc := range missCases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := prepared.Read(tc.path)
			if doc != nil || !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unprepared %q: doc = %v, err = %v", tc.path, doc, err)
			}
			var pathErr *fs.PathError
			if !errors.As(err, &pathErr) || pathErr.Op != "read" || pathErr.Path != tc.path {
				t.Errorf("PathError = %#v, want op=read path=%q", pathErr, tc.path)
			}
		})
	}
	if !slices.Equal(rawCalls, wantCalls) {
		t.Errorf("backing reads after replay and misses = %v, want %v", rawCalls, wantCalls)
	}
}
