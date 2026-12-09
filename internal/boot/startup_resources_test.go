// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func TestStartupEncryptionLog(t *testing.T) {
	for _, tc := range []struct {
		configured, logged string
		mode               int32
	}{
		{"plain", "plaintext", config.EncryptionPlain},
		{"md5", "MD5", config.EncryptionMD5},
		{"SHA1", "SHA1", config.EncryptionSHA1},
		{"sha256", "SHA256", config.EncryptionSHA256},
		{"sha512", "SHA512", config.EncryptionSHA512},
		{"bcrypt", "bcrypt", config.EncryptionPlain},
		{"BcRyPt", "bcrypt", config.EncryptionPlain},
		{"unknown", "plaintext", config.EncryptionPlain},
	} {
		t.Run(tc.configured, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.lua")
			if err := os.WriteFile(path, []byte("encryptionType = '"+tc.configured+"'"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Number(config.Encryption); got != tc.mode {
				t.Fatalf("legacy encryption = %d, want %d", got, tc.mode)
			}
			var out strings.Builder
			s := Server{Config: cfg, out: newConsole(&out)}
			s.logEncryption()
			if want := "> Using " + tc.logged + " encryption\n"; out.String() != want {
				t.Errorf("log = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestLoadConfigInstallsDefaultTemplate(t *testing.T) {
	const template = "sqlType = 'sqlite'\n"
	const existing = "sqlType = 'mysql'\n"
	for _, tc := range []struct {
		name, configFile, existing, want string
		makeTemplate, makeSymlink        bool
	}{
		{name: "copy template", makeTemplate: true, want: template},
		{name: "keep existing", makeTemplate: true, existing: existing, want: existing},
		{name: "keep dangling symlink", makeTemplate: true, makeSymlink: true},
		{name: "explicit default path", makeTemplate: true, configFile: config.DefaultFile},
		{name: "explicit alternate path", makeTemplate: true, configFile: "other.lua"},
		{name: "missing template"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tc.makeTemplate {
				if err := os.WriteFile("config.lua.dist", []byte(template), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.existing != "" {
				if err := os.WriteFile(config.DefaultFile, []byte(tc.existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.makeSymlink {
				if err := os.Symlink("missing.lua", config.DefaultFile); err != nil {
					t.Skipf("cannot create symlink: %v", err)
				}
			}
			var out strings.Builder
			s := &Server{opts: Options{Overrides: config.Overrides{ConfigFile: tc.configFile}}, out: newConsole(&out)}
			// Stop immediately after loading the config, before initializing logs and scripts.
			err := s.loadConfig(&out)
			if err == nil {
				t.Fatal("expected startup to stop without a datapack")
			}
			if tc.want != "" {
				contents, err := os.ReadFile(config.DefaultFile)
				if err != nil || string(contents) != tc.want {
					t.Fatalf("config contents = %q, error = %v, want %q", contents, err, tc.want)
				}
			} else if tc.makeSymlink {
				if target, err := os.Readlink(config.DefaultFile); err != nil || target != "missing.lua" {
					t.Fatalf("config symlink = %q, error = %v", target, err)
				}
			} else if _, err := os.Lstat(config.DefaultFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected missing default config, got %v", err)
			}
			if created := strings.Contains(out.String(), ">> Creating config.lua from config.lua.dist..."); created != (tc.want == template) {
				t.Fatalf("unexpected startup output:\n%s", &out)
			}
		})
	}
}

func TestInstallDefaultConfigRejectsExistingDestination(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("config.lua.dist", []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.DefaultFile, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installDefaultConfig("config.lua.dist", config.DefaultFile); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected exclusive publication to fail, got %v", err)
	}
	if contents, err := os.ReadFile(config.DefaultFile); err != nil || string(contents) != "existing" {
		t.Fatalf("config contents = %q, error = %v", contents, err)
	}
	if temps, err := filepath.Glob(".otz-config-*.tmp"); err != nil || len(temps) != 0 {
		t.Fatalf("temporary config files = %v, error = %v", temps, err)
	}
}

func TestRunfileClosesAfterFailedPIDWrite(t *testing.T) {
	for _, name := range []string{"create", "truncate"} {
		t.Run(name, func(t *testing.T) {
			env := newReservedEnv(t, "")
			dir := filepath.Join(env.dir, "missing")
			path := filepath.Join(dir, "server.pid")
			env.opts.Overrides.RunFile = path

			s := bootTestServer(t, env)
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("Runfile directory should be missing after Boot: %v", err)
			}

			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if name == "truncate" {
				if err := os.WriteFile(path, []byte("1234"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()

			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("runfile after Close: %v", err)
			}
			if len(content) != 0 {
				t.Fatalf("runfile after Close = %q, expected empty", content)
			}
		})
	}
}

func TestRunfileIgnoresShortPath(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "ab"
	const keep = "preservar"
	if err := os.WriteFile("config.lua", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(keep), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadWith("config.lua", config.Overrides{RunFile: path})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Config: cfg}
	s.writeRunfile()
	s.Close()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.runfile != "" || string(content) != keep {
		t.Fatalf("short path: runfile registered = %q, content = %q", s.runfile, content)
	}
}
