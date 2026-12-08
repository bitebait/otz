// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
)

func TestStartupConfigWarnsAboutUTF8InRawMode(t *testing.T) {
	for _, tc := range []struct {
		name, setting, message string
		warn                   bool
	}{
		{"raw UTF-8", "clientEncoding = 'raw'", "Ol\u00e1", true},
		{"default raw UTF-8", "", "Ol\u00e1", true},
		{"conversion enabled", "clientEncoding = 'latin1'", "Ol\u00e1", false},
		{"ASCII", "clientEncoding = 'raw'", "Hello", false},
		{"Latin-1 bytes", "clientEncoding = 'raw'", "Ol\xe1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, fmt.Sprintf("sqlType = 'sqlite'\n%s\nmotd = '%s'\nserverName = '%s'", tc.setting, tc.message, tc.message))
			if err := os.WriteFile("mods/greeting.lua", []byte("print('Ol\u00e1')"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load("entry.lua")
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			s := &Server{out: newConsole(&out)}
			if err := s.checkStartupConfig(cfg); err != nil {
				t.Fatal(err)
			}
			const warning = `> WARNING: "entry.lua" contains non-ASCII UTF-8 text (first at line 3) with clientEncoding = "raw". Set clientEncoding = "latin1" for 8.60 clients that use Latin-1. Run otz --check to inspect text sources.` + "\n"
			var want string
			if tc.warn {
				want = warning
			}
			if out.String() != want {
				t.Fatalf("startup diagnostics = %q, want %q", &out, want)
			}
		})
	}
}

func TestStartupConfigCapsWarnings(t *testing.T) {
	var settings strings.Builder
	settings.WriteString("sqlType = 'SQLite'\nencryptionType = 'typo'\nloginPot = 7171\n")
	for i := range 11 {
		fmt.Fprintf(&settings, "unknownSetting%02d = true\n", i)
	}
	preflightFixture(t, settings.String())
	cfg, err := config.Load("entry.lua")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	s := &Server{out: newConsole(&out)}
	if err := s.checkStartupConfig(cfg); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if strings.Count(text, "> WARNING: ") != 12 || strings.Contains(text, "unknownSetting09") ||
		!strings.Contains(text, "> WARNING: loginPot: unknown configuration key; use loginPort\n") ||
		!strings.Contains(text, "> WARNING: ... and 2 more; run otz --check\n") ||
		!strings.Contains(text, "> WARNING: unknown encryptionType falls back to plain") {
		t.Fatalf("startup diagnostics:\n%s", text)
	}
}

func TestStartupConfigReportsMissingDatapackPaths(t *testing.T) {
	for _, tc := range []struct{ name, path, remedy string }{
		{"data directory", "data", "Set dataDirectory"},
		{"items OTB", "data/items/items.otb", "Install the datapack's items/items.otb"},
		{"items XML", "data/items/items.xml", "Install the datapack's items/items.xml"},
		{"mods directory", "mods", "Create the mods directory"},
		{"map", "data/world/start.otbm", "Set mapName"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preflightFixture(t, "sqlType = 'sqlite'")
			if err := os.RemoveAll(tc.path); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load("entry.lua")
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			s := &Server{out: newConsole(&out)}
			if err := s.checkStartupConfig(cfg); err == nil || !strings.Contains(out.String(), tc.path) || !strings.Contains(out.String(), tc.remedy) {
				t.Fatalf("err = %v, startup diagnostics:\n%s", err, &out)
			}
			s.opts.preparedDatapack = &bootDatapack{}
			if err := s.checkStartupConfig(cfg); err != nil {
				t.Fatalf("startup with a prepared datapack: %v", err)
			}
		})
	}
}
