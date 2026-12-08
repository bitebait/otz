// SPDX-License-Identifier: GPL-3.0-or-later

package datapack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScanEncodingLuaAndXML(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "settings.cfg")
	dataDir := filepath.Join(root, "data")
	modsDir := filepath.Join(root, "mods")
	writeEncodingSource(t, configFile, "\xef\xbb\xbf-- portugu\u00eas\r\nmotd = \"Ol\u00e1 —\"\r\n")
	writeEncodingSource(t, filepath.Join(dataDir, "nested", "strings.LUA"),
		"--[==[\nignored русский\n]==]\n"+
			"local pt = \"Ol\\\"\u00e1\" -- \u00e7\n"+
			"local text = 'Ol\xe1'\n"+
			"local long = [=[\n— “\nł\n]=]\n")
	writeEncodingSource(t, filepath.Join(dataDir, "clean.xml"), "<root text=\"\u00c9t\u00e9&#255;\"/>")
	writeEncodingSource(t, filepath.Join(dataDir, "legacy.lua"), "name = \"Ol\xe1, a\xe7\xe3o\"")
	writeEncodingSource(t, filepath.Join(dataDir, "ignored.txt"), "\"—\"")
	writeEncodingSource(t, filepath.Join(modsDir, "nested", "strings.XML"),
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"+
			"<!-- русский\n— -->\n"+
			"<mod name=\"\u00c9t\u00e9\nł\">\n"+
			"<![CDATA[&#x2014;\n<!-- — -->\n]]>\n"+
			"<text>&#x4E2D; &#8212;</text>\n</mod>")
	result, err := ScanEncoding(configFile, dataDir, modsDir)
	if err != nil {
		t.Fatal(err)
	}
	rel := func(name string) string { return encodingTestPath(t, filepath.Join(root, name)) }
	luaFile := rel("data/nested/strings.LUA")
	xmlFile := rel("mods/nested/strings.XML")
	want := []EncodingFinding{
		{File: luaFile, Line: 4, Rune: 'á', Kind: EncodingLuaUTF8Latin1},
		{File: luaFile, Line: 7, Rune: '—', Kind: EncodingLuaUTF8NonLatin1, HasFallback: true},
		{File: luaFile, Line: 8, Rune: 'ł', Kind: EncodingLuaUTF8NonLatin1},
		{File: xmlFile, Line: 5, Rune: 'ł', Kind: EncodingXMLNonLatin1},
		{File: xmlFile, Line: 7, Rune: '—', Kind: EncodingXMLNonLatin1},
		{File: xmlFile, Line: 9, Rune: '中', Kind: EncodingXMLNonLatin1},
		{File: rel("settings.cfg"), Line: 2, Rune: 'á', Kind: EncodingLuaUTF8Latin1},
	}
	if !slices.Equal(result.Findings, want) || result.Omitted != 0 || len(result.SkippedFiles) != 0 {
		t.Fatalf("scan = %+v, want findings %+v with no omissions", result, want)
	}
}

func TestScanEncodingLuaLiterals(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		runes        []rune
	}{
		{"escaped newline", "local text = \"ASCII\\\r\n\u00e9\"\n", []rune{0, 'é'}},
		{"recover after unterminated short string", "\"broken\nlocal text = '\u00e9'\n", []rune{0, 'é'}},
		{"long comment and literal on same line", "--[=[\u00e9]=] [==[\u00e9]==]\n", []rune{'é'}},
		{"mismatched long delimiters", "[==[\n]=]—\n]==]\n", []rune{0, '—', 0}},
		{"invalid bytes and replacement character", "\"\xff\xef\xbf\xbd\"\n", []rune{0}},
		{"ignore text outside literals", "ł -- ą\nlocal x = [=[中文]=]\n", []rune{0, '中'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lexer luaEncodingLexer
			data := []byte(tc.source)
			for i, want := range tc.runes {
				line, rest := encodingLine(data, true)
				data = rest
				if got := lexer.line(line); got != want {
					t.Errorf("line %d: got %U, want %U", i+1, got, want)
				}
			}
		})
	}
}

func TestScanEncodingXMLCharsets(t *testing.T) {
	for _, tc := range []struct {
		name, label, value string
		want               rune
	}{
		{"Latin-1 literal bytes", "ISO-8859-1", "Ol\xe1\xc5\x82", 0},
		{"Latin-1 alias", "latin1", "\xc5\x82", 0},
		{"ASCII numeric reference", "US-ASCII", "&#8212;", '—'},
		{"Latin-1 numeric reference", "latin-1", "&#x00002014;", '—'},
		{"CP1252 punctuation", "Windows-1252", "\x97", '—'},
		{"CP1252 euro", "cp1252", "\x80", '€'},
		{"Latin-9 ligature", "iso-8859-15", "\xbc", 'Œ'},
		{"Latin-9 unmodified byte", "ISO-8859-15", "\xe9", 0},
		{"UTF-8 Latin-1 text", "UTF-8", "Übergröße", 0},
		{"UTF-8 Cyrillic text", "utf-8", "Русский", 'Р'},
		{"UTF-8 replacement character", "utf-8", "\ufffd", '\ufffd'},
		{"UTF-8 French ligature", "utf-8", "cœur", 'œ'},
		{"invalid numeric references", "ascii", "&#x110000; &#xD800; &#x; &#-1; &#256", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf("<?xml version='1.0' encoding = '%s'?>\n<root value=\"%s\"/>", tc.label, tc.value))
			lexer := xmlEncodingLexer{decode: xmlEncodingDecoder(body)}
			_, line := encodingLine(body, false)
			if got := lexer.line(line); got != tc.want {
				t.Fatalf("scan = %U, want %U", got, tc.want)
			}
		})
	}
}

func TestScanEncodingLimits(t *testing.T) {
	root := t.TempDir()
	for i := range 11 {
		writeEncodingSource(t, filepath.Join(root, fmt.Sprintf("%02d.lua", i)), strings.Repeat("return \"\u00e9 —\"\n", 6))
	}
	bigPath := filepath.Join(root, "large.xml")
	writeEncodingSource(t, bigPath, "")
	if err := os.Truncate(bigPath, maxEncodingFileBytes+1); err != nil {
		t.Fatal(err)
	}
	got, err := ScanEncoding("", root, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Findings) != 50 || got.Omitted != 5 || !slices.Equal(got.SkippedFiles, []string{encodingTestPath(t, bigPath)}) {
		t.Fatalf("got %d findings, %d omitted, and %v skipped", len(got.Findings), got.Omitted, got.SkippedFiles)
	}
	for i, finding := range got.Findings {
		if finding.Line != i%5+1 || finding.Rune != 'é' {
			t.Fatalf("finding %d = %+v, want first character on one of the first five lines", i, finding)
		}
	}
}

func TestScanEncodingGlobalInputLimits(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "script.lua")
	writeEncodingSource(t, path, "return \"\u00e9\"")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		files     int
		bytesLeft int
	}{
		{"byte limit", 0, 5},
		{"file limit", maxEncodingFiles, maxEncodingTotalBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := encodingScan{cwd: cwd, seen: make(map[string]struct{}), bytesLeft: tc.bytesLeft}
			for i := range tc.files {
				scan.seen[fmt.Sprint(i)] = struct{}{}
			}
			if err := scan.file(path, true); err != nil {
				t.Fatal(err)
			}
			if got := scan.result; !slices.Equal(got.SkippedFiles, []string{encodingTestPath(t, path)}) || len(got.Findings) != 0 {
				t.Fatalf("scan beyond input limit = %+v, want skipped file", got)
			}
		})
	}
}

func TestScanEncodingRetainsResultsAfterReadError(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing.lua")
	good := filepath.Join(root, "script.lua")
	writeEncodingSource(t, good, "return \"—\"")
	got, err := ScanEncoding(missing, root, "")
	want := []EncodingFinding{{File: encodingTestPath(t, good), Line: 1, Rune: '—', Kind: EncodingLuaUTF8NonLatin1, HasFallback: true}}
	if !errors.Is(err, fs.ErrNotExist) || !slices.Equal(got.Findings, want) {
		t.Fatalf("scan = %+v, %v, want %+v and an error for the missing file", got, err, want)
	}
}

func writeEncodingSource(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func encodingTestPath(t *testing.T, path string) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}
