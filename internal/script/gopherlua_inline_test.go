// SPDX-License-Identifier: GPL-3.0-or-later

package script

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGopherLuaInlineConsistency(t *testing.T) {
	python := python3Path(t.Context())
	if python == "" {
		t.Skip("Python 3.7 or later is required to run go-inline")
	}
	gofmt, err := exec.LookPath("gofmt")
	if err != nil {
		t.Skip("gofmt is required to compare go-inline output")
	}
	// Capture generator writes in memory so the vendored sources are read-only.
	const check = `
from contextlib import nullcontext
from glob import glob
from io import StringIO
from pathlib import Path
import subprocess
import sys

def capture_open(name, mode="r"):
    if mode == "w":
        generated[name] = StringIO()
        return nullcontext(generated[name])
    return open(name, mode)

gofmt = sys.argv[1]
sys.argv = ["./_tools/go-inline", *sorted(glob("*.go"))]
generated = {}
exec(compile(Path(sys.argv[0]).read_bytes(), sys.argv[0], "exec"), {"open": capture_open})
for name in ("state.go", "vm.go"):
    source = generated[name].getvalue().encode()
    formatted = subprocess.run([gofmt], input=source, stdout=subprocess.PIPE, check=True).stdout
    if formatted != Path(name).read_bytes().replace(b"\r\n", b"\n"):
        sys.exit(name + " differs from go-inline output")
`
	cmd := exec.CommandContext(t.Context(), python, "-I", "-W", "ignore::SyntaxWarning", "-c", check, gofmt)
	cmd.Dir = filepath.Join("..", "..", "third_party", "gopher-lua")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go-inline consistency: %v\n%s", err, out)
	}
}

func python3Path(ctx context.Context) string {
	return resolvePython3(func(name string) (string, []byte, error) {
		cmd := exec.CommandContext(ctx, name, "-I", "-c", "import sys; print(sys.version_info[0] if sys.version_info >= (3, 7) else 0)")
		out, err := cmd.Output()
		return cmd.Path, out, err
	})
}

func resolvePython3(probe func(string) (string, []byte, error)) string {
	for _, name := range []string{"python3", "python"} {
		path, version, err := probe(name)
		if err == nil && strings.TrimSpace(string(version)) == "3" {
			return path
		}
	}
	return ""
}

func TestResolvePython3(t *testing.T) {
	for _, tc := range []struct {
		name, first, fallback, want string
	}{
		{"missing executables", "missing", "missing", ""},
		{"store launcher fails", "stub", "missing", ""},
		{"python 2 is rejected", "missing", "2", ""},
		{"fallback after an older python 3", "0", "3", "bin/python"},
		{"silent launcher is rejected", "", "missing", ""},
		{"python3 is preferred", "3", "3", "bin/python3"},
		{"python alias is accepted", "missing", "3", "bin/python"},
		{"fallback after store launcher", "stub", "3", "bin/python"},
		{"fallback after python 2", "2", "3", "bin/python"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolvePython3(func(name string) (string, []byte, error) {
				version := tc.first
				if name == "python" {
					version = tc.fallback
				}
				switch version {
				case "missing":
					return "", nil, exec.ErrNotFound
				case "stub":
					return "bin/" + name, nil, errors.New("launcher failed")
				}
				return "bin/" + name, []byte(version + "\r\n"), nil
			})
			if got != tc.want {
				t.Fatalf("resolved interpreter = %q, want %q", got, tc.want)
			}
		})
	}
}
