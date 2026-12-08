// SPDX-License-Identifier: GPL-3.0-or-later

package boot

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/bitebait/otz/internal/config"
	"github.com/bitebait/otz/internal/textlog"
)

func TestBannerLayout(t *testing.T) {
	for _, tc := range []struct {
		name, version, toolchain string
		settings                 []debug.BuildSetting
		want                     string
	}{
		{"clean revision", "0.1.0", "go1.27", []debug.BuildSetting{{Key: "vcs.revision", Value: "0453cf8c1234"}}, "OTZ 0.1.0 (0453cf8, go1.27)"},
		{"dirty revision", "0.1.0", "go1.27", []debug.BuildSetting{{Key: "vcs.revision", Value: "0453cf8c1234"}, {Key: "vcs.modified", Value: "true"}}, "OTZ 0.1.0 (0453cf8-dirty, go1.27)"},
		{"unavailable revision", "0.1.0", "go1.27", nil, "OTZ 0.1.0 (go1.27)"},
		{"dirty without revision", "0.1.0", "go1.27", []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}, "OTZ 0.1.0 (go1.27)"},
		{"empty revision", "0.1.0", "go1.27", []debug.BuildSetting{{Key: "vcs.revision"}}, "OTZ 0.1.0 (go1.27)"},
		{"custom build", strings.Repeat("a", 80), "devel \u2603\x1b" + strings.Repeat("b", 80), nil, "OTZ aaaaa... (devel ??" + strings.Repeat("b", 19) + "...)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			banner := renderBanner(tc.version, tc.toolchain, tc.settings)
			for i, b := range []byte(banner) {
				if b != '\n' && (b < ' ' || b > '~') {
					t.Fatalf("byte %d is outside printable ASCII: %q", i, b)
				}
			}
			lines := strings.Split(strings.TrimSuffix(banner, "\n"), "\n")
			if len(lines) != 6 || lines[0] != "   ___   _____   _____" {
				t.Fatalf("banner has unexpected layout:\n%s", banner)
			}
			width := 64
			for i, want := range []string{
				tc.want,
				"Protocol 8.60 (TFS 0.4) | " + runtime.GOOS + "/" + runtime.GOARCH,
				"By BiteBait & OTZ Contributors",
				"GPL-3.0 | github.com/bitebait/otz",
			} {
				line := lines[i+1]
				if len(line) < 27 || len(line) > 72 || line[24:] != "|  "+want {
					t.Errorf("line %d = %q, want %q starting at column 25", i+2, line, "|  "+want)
				}
				width = max(width, len(line))
			}
			if lines[5] != strings.Repeat("-", width) {
				t.Errorf("separator = %q, want %d dashes", lines[5], width)
			}
		})
	}
}

func TestBannerConsoleColors(t *testing.T) {
	const cyan, gray, reset = "\x1b[36m", "\x1b[90m", "\x1b[0m"
	banner := startupBanner()
	plain := strings.Split(banner, "\n")
	var console bytes.Buffer
	separator := strings.Repeat("-", 64) + "\n"
	if _, err := io.WriteString(ansiOutput{&console}, banner+separator); err != nil {
		t.Fatal(err)
	}
	colored := strings.Split(console.String(), "\n")
	if colored[0] != cyan+plain[0]+reset {
		t.Errorf("top row = %q", colored[0])
	}
	for i := 1; i < 5; i++ {
		want := cyan + plain[i][:24] + reset + gray + "|" + reset + plain[i][25:]
		if colored[i] != want {
			t.Errorf("row %d = %q, want %q", i+1, colored[i], want)
		}
	}
	if colored[5] != gray+plain[5]+reset || colored[6]+"\n" != separator {
		t.Errorf("separators = %q and %q", colored[5], colored[6])
	}

	console.Reset()
	out, restore := cliOutput(&console, false)
	t.Cleanup(restore)
	if _, err := io.WriteString(out, banner); err != nil {
		t.Fatal(err)
	}
	if console.String() != banner {
		t.Errorf("redirected banner = %q", console.String())
	}

	console.Reset()
	s, err := Boot(Options{
		Overrides: config.Overrides{ConfigFile: filepath.Join(t.TempDir(), "missing.lua")},
		Stdin:     strings.NewReader("y\n"),
		Stdout:    ansiOutput{&console},
	})
	if err == nil {
		s.Close()
		t.Fatal("boot succeeded with a missing config")
	}
	if !strings.Contains(console.String(), strings.Join(colored[:6], "\n")+"\n\n") {
		t.Errorf("startup did not write the colored banner as one block: %q", console.String())
	}
}

func TestStartupWithoutColor(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "stdout.txt")
	out, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	missing := filepath.Join(t.TempDir(), "missing.lua")
	if code := Main([]string{"--no-color", "--config=" + missing}, strings.NewReader("y\n"), out); code != 1 {
		t.Fatalf("exit code = %d, want 1 for missing config", code)
	}
	got, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.ContainsRune(got, '\x1b') || !bytes.Contains(got, []byte(startupBanner())) {
		t.Errorf("startup console = %q", got)
	}
}

func TestOutputLogStaysPlainWithConsoleColors(t *testing.T) {
	var console bytes.Buffer
	dir := t.TempDir()
	logger := textlog.New(textlog.Options{LogsDir: dir + string(os.PathSeparator), OutputLog: "output.log", ConfigLoaded: true, Console: ansiOutput{&console}})
	if err := logger.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.Close)
	banner := startupBanner()
	logger.Printf("%sWARN sample\n", banner)
	logger.Close()
	logged, err := os.ReadFile(filepath.Join(dir, "output.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(console.String(), "\x1b[33mWARN \x1b[0msample") || bytes.ContainsRune(logged, '\x1b') {
		t.Errorf("console = %q, log = %q", console.String(), logged)
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(banner, "\n")+"\nWARN sample", "\n") {
		if !bytes.Contains(logged, []byte("] "+line+"\n")) {
			t.Errorf("log is missing %q", line)
		}
	}
}
