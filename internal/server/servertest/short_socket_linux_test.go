//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package servertest

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortSocketDirUsesTheEnvironmentWhenItFits(t *testing.T) {
	// The process temporary directory can be longer than a pathname socket.
	// A short unique directory still fits, and two runs do not share it.
	t.Setenv("GOTMPDIR", "/tmp")
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)

	first := ShortSocketDir(t)
	second := ShortSocketDir(t)
	if first == second {
		t.Fatalf("directories are not unique: %s", first)
	}
	for _, dir := range []string{first, second} {
		rel, err := filepath.Rel(parent, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			t.Fatalf("dir = %s, want a child of %s", dir, parent)
		}
		if !strings.HasPrefix(filepath.Base(dir), "o") {
			t.Fatalf("name = %s, want prefix o", filepath.Base(dir))
		}
		fi, err := os.Lstat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("mode = %o, want 0700", fi.Mode().Perm())
		}
		if got := len(filepath.Join(dir, unixSocketFile)); got > unixPathMax {
			t.Fatalf("socket path length = %d", got)
		}
	}
}

func TestShortSocketDirFallsBackWhenTheEnvironmentIsTooLong(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("e", 90))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)

	dir := ShortSocketDir(t)
	rel, err := filepath.Rel(long, dir)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		t.Fatalf("long temp was used: %s", dir)
	}
	entries, err := os.ReadDir(long)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("long candidate left behind: %d", len(entries))
	}
	if got := len(filepath.Join(dir, unixSocketFile)); got > unixPathMax {
		t.Fatalf("socket path length = %d", got)
	}
}

func TestShortSocketDirAcceptsAPathnameSocket(t *testing.T) {
	dir := ShortSocketDir(t)
	path := filepath.Join(dir, unixSocketFile)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	_ = c.Close()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestShortSocketDirRemovesTheDirectory(t *testing.T) {
	var dir string
	t.Run("create", func(t *testing.T) {
		dir = ShortSocketDir(t)
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory %s after cleanup: %v", dir, err)
	}
}
