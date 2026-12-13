//go:build linux

// SPDX-License-Identifier: GPL-3.0-or-later

package servertest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// unixPathMax is the pathname capacity of sockaddr_un on Linux, excluding the NUL.
const unixPathMax = 107

// unixSocketFile is the longest final component callers append under the directory.
const unixSocketFile = "control.sock"

// ShortSocketDir creates a mode 0700 directory for a pathname Unix socket and
// removes it when the test ends. The process temporary directory is used when
// a socket named control.sock still fits. A shorter directory is used when it
// does not.
func ShortSocketDir(t *testing.T) string {
	t.Helper()
	var last error
	for _, parent := range socketParents() {
		// "o" keeps the directory name short enough for sockaddr_un.
		// MkdirTemp makes the name unique without a shared counter.
		dir, err := os.MkdirTemp(parent, "o")
		if err != nil {
			last = err
			continue
		}
		if len(filepath.Join(dir, unixSocketFile)) > unixPathMax {
			if err := os.RemoveAll(dir); err != nil {
				last = err
			} else {
				last = errors.New("path does not fit in sockaddr_un")
			}
			continue
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	if last == nil {
		last = errors.New("path does not fit in sockaddr_un")
	}
	t.Fatalf("unix socket directory: %v", last)
	return ""
}

func socketParents() []string {
	var out []string
	seen := make(map[string]struct{})
	for _, parent := range []string{os.TempDir(), "/tmp", "/var/tmp"} {
		parent = filepath.Clean(parent)
		if parent == "." {
			continue
		}
		if _, ok := seen[parent]; ok {
			continue
		}
		seen[parent] = struct{}{}
		out = append(out, parent)
	}
	return out
}
