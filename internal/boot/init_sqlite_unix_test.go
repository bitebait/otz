// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || darwin

package boot

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameSQLiteExclusive(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source.sqlite"), filepath.Join(dir, "new.sqlite")
	if err := os.WriteFile(src, []byte("database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameSQLiteExclusive(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source after rename: %v", err)
	}
	if err := os.WriteFile(src, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameSQLiteExclusive(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing destination: %v", err)
	}
	if contents, err := os.ReadFile(src); err != nil || string(contents) != "replacement" {
		t.Fatalf("source contents after refusal = %q, err = %v", contents, err)
	}
	if contents, err := os.ReadFile(dst); err != nil || string(contents) != "database" {
		t.Fatalf("destination contents = %q, err = %v", contents, err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("destination permissions = %o", info.Mode().Perm())
	}
}
