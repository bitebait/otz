// SPDX-License-Identifier: GPL-3.0-or-later

package luavm

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadDataDirectoryConfiguredPrefix(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "packs", "Custom")
	for _, dir := range []string{
		"packs/Custom", "packs/Custom/probe", "packs/Custom_x/probe",
		"packs/Custom/packs/Custom_x/probe", "outside",
	} {
		dir = filepath.FromSlash(dir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "marker.lua"), []byte("entered = true"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name, root, dir string
		want            bool
	}{
		{"absolute root", data, data, true},
		{"absolute prefix", data, data + "//probe/", true},
		{"repeated separators", data, base + "//packs//Custom//probe/", true},
		{"case of the prefix", data, strings.ToUpper(data) + "/probe/", runtime.GOOS == "windows"},
		{"relative prefix", "packs/Custom/", "./packs//Custom/probe/", true},
		{"relative to data", data, "probe/", true},
		{"legacy prefix", data, "data/probe/", true},
		{"absolute partial prefix", data, data + "_x/probe/", false},
		{"relative partial prefix", "packs/Custom/", "packs/Custom_x/probe/", false},
		{"outside", data, filepath.Join(base, "outside"), false},
		{"parent before cleaning", data, data + "/probe/../probe/", false},
		{"colon", data, data + "/probe:other/", false},
		{"nul", data, data + "/probe\x00/", false},
	}
	in, _ := newTestInterface(t, "")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !in.LoadBuffer("entered = false") {
				t.Fatal("could not reset the marker")
			}
			loaded := in.LoadDataDirectory(tt.root, tt.dir, false)
			if entered := in.GlobalBool("entered", false); loaded != tt.want || entered != tt.want {
				t.Errorf("loaded = %t, entered = %t, want both %t", loaded, entered, tt.want)
			}
		})
	}
}

func TestLoadDataDirectoryRejectsLinks(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "pack")
	for _, dir := range []string{"pack/real/child", "pack/nested/sub", "pack/internal", "pack/external", "pack/boot", "outside"} {
		if err := os.MkdirAll(filepath.Join(base, filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"pack/real/child/marker.lua", "outside/marker.lua"} {
		if err := os.WriteFile(filepath.Join(base, filepath.FromSlash(name)), []byte("entered = true"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "real", "x.lua"), []byte("rootLoaded = true"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, link := range [][2]string{
		{"pack/real", "root-link"},
		{"pack/real", "pack/alias"},
		{"outside", "pack/nested/sub/alias"},
		{"pack/real/child/marker.lua", "pack/internal/marker.lua"},
		{"outside/marker.lua", "pack/external/marker.lua"},
		{"pack/real/child/marker.lua", "pack/boot/marker.lua"},
		{"pack/real/child", "pack/boot/directory.lua"},
	} {
		err := os.Symlink(filepath.Join(base, filepath.FromSlash(link[0])), filepath.Join(base, filepath.FromSlash(link[1])))
		if err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("creating links requires Windows Developer Mode or privileges: %v", err)
			}
			t.Fatal(err)
		}
	}

	in, _ := newTestInterface(t, "")
	if !in.LoadDataDirectory(data, "nested", false) {
		t.Fatal("nonrecursive loading examined a nested link")
	}
	for _, tt := range []struct{ root, dir string }{
		{data, "alias/child"},
		{data, filepath.Join(data, "alias", "child")},
		{data, "nested"},
		{data, "internal"},
		{data, "external"},
	} {
		if in.LoadDataDirectory(tt.root, tt.dir, true) || in.GlobalBool("entered", false) {
			t.Errorf("followed a link loading %q relative to %q", tt.dir, tt.root)
		}
	}
	rootLink := filepath.Join(base, "root-link") + string(os.PathSeparator)
	if !in.LoadDataDirectory(rootLink, ".", false) || !in.GlobalBool("rootLoaded", false) {
		t.Fatal("loading through the configured root link did not execute x.lua")
	}
	if !in.LoadDataDirectory(rootLink, rootLink+"child/", false) || !in.GlobalBool("entered", false) {
		t.Fatal("the configured root prefix did not resolve through the root link")
	}
	if !in.LoadDataDirectory(data, "data/real/child", false) || !in.GlobalBool("entered", false) {
		t.Fatal("data prefix did not resolve relative to the configured directory")
	}
	boot, _ := newTestInterface(t, "")
	if !boot.LoadDirectory(filepath.Join(data, "boot")) || !boot.GlobalBool("entered", false) {
		t.Fatal("boot loading did not follow the file link and skip the directory link")
	}
}
