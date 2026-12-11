// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportBoundaries(t *testing.T) {
	const module = "example.org/engine"
	worldFile := filepath.Join("internal", "world", "world.go")
	tilesFile := filepath.Join("internal", "world", "mapdata", "tiles.go")
	windowsFile := filepath.Join("internal", "netmsg", "wire_windows.go")
	brokenFile := filepath.Join("internal", "position", "broken.go")
	cases := []struct {
		name, file, source, diagnostic string
		status                         int
	}{
		{name: "standard library", file: worldFile, source: "package world\nimport \"net\"\n"},
		{name: "similar package", file: worldFile, source: "package world\nimport \"" + module + "/internal/netmsg\"\n"},
		{name: "other module", file: worldFile, source: "package world\nimport \"example.org/other/internal/db\"\n"},
		{name: "exact import", file: worldFile, source: "package world\nimport \"" + module + "/internal/db\"\n",
			diagnostic: filepath.ToSlash(worldFile) + ":2:8: prohibited import", status: 1},
		{name: "alias in subpackage", file: tilesFile, source: "package mapdata\nimport sockets \"" + module + "/internal/net/tcp\"\n",
			diagnostic: filepath.ToSlash(tilesFile) + ":2:16: prohibited import", status: 1},
		{name: "blank import on Windows", file: windowsFile,
			source:     "//go:build windows\n\npackage netmsg\nimport _ \"" + module + "/internal/server\"\n",
			diagnostic: filepath.ToSlash(windowsFile) + ":4:10: prohibited import", status: 1},
		{name: "test file", file: filepath.Join("internal", "world", "world_test.go"), source: "package world\nimport \"" + module + "/internal/db\"\n"},
		{name: "testdata directory", file: filepath.Join("internal", "world", "testdata", "example.go"), source: "invalid Go"},
		{name: "invalid import syntax", file: brokenFile, source: "package position\nimport (\n",
			diagnostic: filepath.ToSlash(brokenFile) + ":2:", status: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, "go.mod", "module \""+module+"\" // local module\n\n")
			for _, dir := range []string{"world", "netmsg", "position"} {
				if err := os.MkdirAll(filepath.Join(root, "internal", dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			writeFixture(t, root, tc.file, tc.source)
			var out bytes.Buffer
			if status := run(root, &out); status != tc.status {
				t.Fatalf("status = %d, want %d; diagnostics: %s", status, tc.status, &out)
			}
			if tc.diagnostic == "" && out.Len() != 0 || !strings.Contains(out.String(), tc.diagnostic) {
				t.Errorf("diagnostics = %q, want %q", &out, tc.diagnostic)
			}
		})
	}
}

func TestImportLintRejectsInvalidRoot(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if status := run(root, &out); status != 2 || !strings.Contains(out.String(), "go.mod") {
		t.Fatalf("status = %d, diagnostics: %s", status, &out)
	}
}

func writeFixture(t *testing.T, root, path, contents string) {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}
